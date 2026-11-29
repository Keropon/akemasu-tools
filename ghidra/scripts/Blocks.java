// Blocks.java - list memory blocks (name, start, end, size).
import ghidra.app.script.GhidraScript;
import ghidra.program.model.listing.*;
import ghidra.program.model.mem.*;

public class Blocks extends GhidraScript {
    public void run() throws Exception {
        for (MemoryBlock blk : currentProgram.getMemory().getBlocks()) {
            println(blk.getName() + "  " + blk.getStart() + "  " + blk.getEnd() + "  size=" + blk.getSize() + "  r=" + blk.isRead() + " w=" + blk.isWrite() + " x=" + blk.isExecute());
        }
        println("imagebase=" + currentProgram.getImageBase());
    }
}